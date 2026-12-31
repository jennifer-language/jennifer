// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

// Responses the program sends in parts (httpd.respondStream) and connections it
// takes over (httpd.upgrade).
//
// The ResponseWriter stays with the handler goroutine here too: httpd.write,
// flush and close hand it their work over streamState.ops and wait for the
// result. Only the write deadline is set from elsewhere, which net/http allows,
// to end a write that is blocked.

package httpdlib

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	netlib "jennifer-lang.dev/jennifer/internal/lib/net"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// defaultMaxStreams caps the streaming responses and upgraded connections of
// one server (httpd.Options.maxStreams overrides it). They hold no in-flight
// slot, so without a cap clients could open them until descriptors run out.
const defaultMaxStreams = 256

// streamPiece is how much of one httpd.write goes out under one idle timeout:
// a client that takes a large write slowly but steadily is not cut off.
const streamPiece = 32 << 10

// maxEndedStreams bounds the record of how streams ended (endedStreams).
const maxEndedStreams = 4096

type streamOpKind int

const (
	opWrite streamOpKind = iota
	opFlush
	opClose
)

// streamOp is one call's work for the handler goroutine; done receives its
// result.
type streamOp struct {
	kind streamOpKind
	data []byte
	done chan error
}

// streamEnd is why a stream ended other than by httpd.close.
type streamEnd struct {
	kind, msg string
	// told is set once a call has thrown it, so the close that cleans up after
	// that is quiet.
	told bool
}

func (e *streamEnd) err(fnName string) error {
	return runtime.KindedError(e.kind, fnName+": "+e.msg)
}

// streamState is one streaming response.
type streamState struct {
	id      int64
	rs      *reqState
	started chan error // the head's result, for respondStream
	ops     chan streamOp
	stop    chan struct{} // closed by cut
	ended   chan struct{} // closed once the handler takes no more ops

	// length is the Content-Length the program declared, -1 without one (or
	// for a HEAD answer, whose body is never sent); sent counts against it.
	// Both belong to the handler goroutine.
	length, sent int64

	mu   sync.Mutex
	over bool       // the handler is done: rc must not be touched any more
	end  *streamEnd // the reason, when cut or failed
	rc   *http.ResponseController
	idle time.Duration // bounds each piece of a write; 0 none
	// deadline ends the whole stream when it fires (httpd.setWriteDeadline).
	deadline *time.Timer
}

var (
	streamsMu    sync.Mutex
	streams      = map[int64]*streamState{}
	nextStreamID int64
	// endedStreams remembers (boundedly, oldest first out) why a stream ended
	// other than by httpd.close, so its next call says so.
	endedStreams     = map[int64]*streamEnd{}
	endedStreamOrder []int64
)

func resetStreams() {
	streamsMu.Lock()
	defer streamsMu.Unlock()
	streams = map[int64]*streamState{}
	nextStreamID = 0
	endedStreams = map[int64]*streamEnd{}
	endedStreamOrder = nil
}

// resolveCount applies the caps' rules to an httpd.Options field that counts
// something: 0 is def and math.MAX_INT is no limit.
func resolveCount(name string, n, def int64) (int64, error) {
	if n < 0 {
		return 0, fmt.Errorf("%s must be >= 0 (0 selects the default %d, %d = none), got %d", name, def, int64(math.MaxInt64), n)
	}
	if n == 0 {
		return def, nil
	}
	return n, nil
}

// takeStream takes one of the server's maxStreams places, or fails with kind
// "limit".
func (st *serverState) takeStream(fnName string) error {
	for {
		cur := st.streams.Load()
		if cur >= st.maxStreams {
			return limits.Capf("%s: the server already has %d open streams and upgraded connections (httpd.Options.maxStreams)", fnName, st.maxStreams)
		}
		if st.streams.CompareAndSwap(cur, cur+1) {
			return nil
		}
	}
}

func (st *serverState) freeStream() { st.streams.Add(-1) }

// claim marks the request as answered by a stream or an upgrade, after taking a
// place for it. set stores what the handler goroutine is to do. The caller must
// not hold rs.mu.
func (rs *reqState) claim(fnName string, set func()) error {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if rs.responded {
		return answeredErr(fnName, rs)
	}
	if err := rs.srv.takeStream(fnName); err != nil {
		return err
	}
	rs.responded = true
	set()
	close(rs.done)
	return nil
}

// takeHeadersArg reads the `map of string to string` of respondStream and
// upgrade, under setHeader's rules.
func takeHeadersArg(fnName string, v Value) ([]respHeader, error) {
	if v.Kind != runtime.KindMap {
		return nil, fmt.Errorf("%s: headers must be map of string to string, got %s", fnName, v.Kind)
	}
	var out []respHeader
	for _, e := range v.Map() {
		if e.Key.Kind != runtime.KindString || e.Value.Kind != runtime.KindString {
			return nil, fmt.Errorf("%s: headers must be map of string to string, got a %s to %s entry", fnName, e.Key.Kind, e.Value.Kind)
		}
		h := respHeader{key: e.Key.Str(), value: e.Value.Str()}
		if err := checkRespHeader(fnName, h.key, h.value); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, nil
}

// answerArgs reads the arguments respondStream and upgrade share.
func answerArgs(fnName string, args []Value) (*reqState, int64, []respHeader, error) {
	if len(args) != 3 {
		return nil, 0, nil, fmt.Errorf("%s expects 3 arguments (httpd.Request, status, headers), got %d", fnName, len(args))
	}
	rs, err := reqField(fnName, args)
	if err != nil {
		return nil, 0, nil, err
	}
	status, err := takeIntArg(fnName, args, 1, "status")
	if err != nil {
		return nil, 0, nil, err
	}
	headers, err := takeHeadersArg(fnName, args[2])
	if err != nil {
		return nil, 0, nil, err
	}
	return rs, status, headers, nil
}

// lastHeader is the value a client sees of a header set possibly more than once
// (applyHeaders), "" when it is not set.
func lastHeader(headers []respHeader, name string) (string, bool) {
	for i := len(headers) - 1; i >= 0; i-- {
		if strings.EqualFold(headers[i].key, name) {
			return headers[i].value, true
		}
	}
	return "", false
}

// -------- streaming --------

// respondStreamFn implements `httpd.respondStream(req, status, headers) ->
// httpd.Stream`: it sends the response head, with the headers set so far and
// then the given ones, and returns the stream its body is written to.
func respondStreamFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "httpd.respondStream"
	rs, status, headers, err := answerArgs(fn, args)
	if err != nil {
		return runtime.Null(), err
	}
	if status < 200 || status > 999 {
		return runtime.Null(), fmt.Errorf("%s: status %d out of range [200, 999] (a 1xx is not a final response; httpd.upgrade sends a 101)", fn, status)
	}
	if status == http.StatusNoContent || status == http.StatusNotModified {
		return runtime.Null(), fmt.Errorf("%s: a %d response has no body to stream; use httpd.respond", fn, status)
	}
	s := &streamState{
		rs:      rs,
		started: make(chan error, 1),
		ops:     make(chan streamOp),
		stop:    make(chan struct{}),
		ended:   make(chan struct{}),
		length:  -1,
		idle:    rs.srv.writeTimeout,
	}
	rs.mu.Lock()
	declared, ok := lastHeader(append(append([]respHeader(nil), rs.respHeaders...), headers...), "Content-Length")
	rs.mu.Unlock()
	if ok {
		n, err := strconv.ParseUint(declared, 10, 63)
		if err != nil {
			return runtime.Null(), fmt.Errorf("%s: the Content-Length header %q is not a length", fn, declared)
		}
		if rs.r.Method != http.MethodHead {
			s.length = int64(n)
		}
	}
	err = rs.claim(fn, func() {
		rs.status = int(status)
		rs.respHeaders = append(rs.respHeaders, headers...)
		rs.stream = s
	})
	if err != nil {
		return runtime.Null(), err
	}
	// Bounded by the head's write timeout.
	if err := <-s.started; err != nil {
		return runtime.Null(), err
	}
	return makeStream(s.id), nil
}

// serveStream runs a streaming response on the handler goroutine: it sends the
// head, gives the in-flight slot back and then does what the program asks until
// the stream ends. A stream that does not end with httpd.close panics with
// http.ErrAbortHandler, so the client sees a broken transfer and not a short
// response that looks complete.
func (st *serverState) serveStream(w http.ResponseWriter, r *http.Request, rc *http.ResponseController, s *streamState, status int, releaseSlot func()) {
	defer st.freeStream()
	s.mu.Lock()
	s.rc = rc
	s.mu.Unlock()

	_ = rc.SetWriteDeadline(time.Now().Add(st.writeTimeout))
	w.WriteHeader(status)
	if err := rc.Flush(); err != nil {
		s.fail(st, err)
		s.finish()
		s.started <- s.end.err("httpd.respondStream")
		panic(http.ErrAbortHandler)
	}
	_ = rc.SetWriteDeadline(time.Time{})
	releaseSlot()

	streamsMu.Lock()
	nextStreamID++
	s.id = nextStreamID
	streams[s.id] = s
	streamsMu.Unlock()
	s.started <- nil

	closed := false
	defer func() {
		s.finish()
		if !closed {
			panic(http.ErrAbortHandler)
		}
		// net/http still has to write the end of the body.
		_ = rc.SetWriteDeadline(time.Now().Add(st.writeTimeout))
	}()
	for {
		select {
		case <-st.killed:
			s.cut("closed", "the server was shut down")
			return
		case <-s.stop:
			return
		case <-r.Context().Done():
			s.cut("closed", "the client closed the connection")
			return
		case op := <-s.ops:
			err := s.run(st, w, r, op)
			closed = op.kind == opClose && err == nil
			if closed || s.isCut() {
				s.finish() // before the caller goes on, so its next call sees it
				op.done <- err
				return
			}
			op.done <- err
		}
	}
}

// run does one op on the handler goroutine. An error that ends the stream
// leaves it cut.
func (s *streamState) run(st *serverState, w http.ResponseWriter, r *http.Request, op streamOp) error {
	if r.Context().Err() != nil {
		s.cut("closed", "the client closed the connection")
	}
	if s.isCut() {
		return s.tell(op.fn())
	}
	defer s.arm(false)
	switch op.kind {
	case opWrite:
		if s.length >= 0 && int64(len(op.data)) > s.length-s.sent {
			return fmt.Errorf("httpd.write: %d more bytes would pass the Content-Length of %d (%d sent)", len(op.data), s.length, s.sent)
		}
		for data := op.data; len(data) > 0; {
			piece := data[:min(len(data), streamPiece)]
			s.arm(true)
			n, err := w.Write(piece)
			s.sent += int64(n)
			if err != nil {
				s.fail(st, err)
				return s.tell(op.fn())
			}
			data = data[len(piece):]
		}
		return nil
	case opClose:
		if s.length >= 0 && s.sent < s.length {
			s.cut("closed", "the response was cut off short of its Content-Length")
			s.told()
			return fmt.Errorf("httpd.close: the Content-Length is %d, but only %d bytes were written; the connection is closed", s.length, s.sent)
		}
	}
	s.arm(true)
	if err := http.NewResponseController(w).Flush(); err != nil {
		s.fail(st, err)
	}
	if s.isCut() { // also by a deadline that passed meanwhile
		return s.tell(op.fn())
	}
	return nil
}

func (op streamOp) fn() string {
	return [...]string{opWrite: "httpd.write", opFlush: "httpd.flush", opClose: "httpd.close"}[op.kind]
}

// arm sets the write deadline for one piece from the idle timeout, or clears it
// after an op: over HTTP/2 an expired one resets a stream that is only quiet.
// A cut stream keeps the deadline cut has set.
func (s *streamState) arm(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.over || s.end != nil {
		return
	}
	var when time.Time
	if on && s.idle > 0 {
		when = time.Now().Add(s.idle)
	}
	_ = s.rc.SetWriteDeadline(when)
}

// cut ends the stream for the given reason, waking a write that is blocked. The
// first reason stays.
func (s *streamState) cut(kind, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.over || s.end != nil {
		return
	}
	s.end = &streamEnd{kind: kind, msg: msg}
	close(s.stop)
	_ = s.rc.SetWriteDeadline(time.Unix(1, 0))
}

func (s *streamState) isCut() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.end != nil
}

// fail cuts the stream after a failed write: over a deadline that is "timeout",
// anything else means there is no client any more.
func (s *streamState) fail(st *serverState, err error) {
	select {
	case <-st.killed:
		s.cut("closed", "the server was shut down")
		return
	default:
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		s.cut("timeout", "write timed out: the client stopped reading")
		return
	}
	s.cut("closed", "the client closed the connection")
}

// tell is the error of a cut stream for the call fnName.
func (s *streamState) tell(fnName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.end.told = true
	return s.end.err(fnName)
}

func (s *streamState) told() {
	s.mu.Lock()
	s.end.told = true
	s.mu.Unlock()
}

// finish retires the stream: from here on nothing touches the connection, which
// may already serve its next request. A second call does nothing.
func (s *streamState) finish() {
	s.mu.Lock()
	if s.over {
		s.mu.Unlock()
		return
	}
	s.over = true
	if s.deadline != nil {
		s.deadline.Stop()
	}
	end := s.end
	s.mu.Unlock()
	streamsMu.Lock()
	delete(streams, s.id)
	if end != nil && s.id != 0 {
		endedStreams[s.id] = end
		endedStreamOrder = append(endedStreamOrder, s.id)
		if len(endedStreamOrder) > maxEndedStreams {
			delete(endedStreams, endedStreamOrder[0])
			endedStreamOrder = endedStreamOrder[1:]
		}
	}
	streamsMu.Unlock()
	close(s.ended)
}

// endedErr is the error of a call on a stream that is not open: why it ended,
// or that the program closed it.
func endedErr(fnName string, id int64) error {
	if id == 0 {
		return fmt.Errorf("%s: httpd.Stream is unset (a zero value, not one httpd.respondStream returned)", fnName)
	}
	streamsMu.Lock()
	defer streamsMu.Unlock()
	if end := endedStreams[id]; end != nil {
		end.told = true
		return end.err(fnName)
	}
	return runtime.KindedError("closed", fmt.Sprintf("%s: httpd.Stream id %d is not open (already closed)", fnName, id))
}

// openStream resolves a call's httpd.Stream argument.
func openStream(fnName string, v Value) (*streamState, int64, error) {
	id, err := extractID(fnName, "Stream", v)
	if err != nil {
		return nil, 0, err
	}
	streamsMu.Lock()
	s := streams[id]
	streamsMu.Unlock()
	if s == nil {
		return nil, id, endedErr(fnName, id)
	}
	return s, id, nil
}

// errStreamEnded is do's result when the stream ended before it took the op,
// after the caller had looked it up.
var errStreamEnded = errors.New("the stream has ended")

// send is do for write and flush, for which an ended stream is an error.
func (s *streamState) send(op streamOp, cancel <-chan struct{}) error {
	err := s.do(op, cancel)
	if err == errStreamEnded {
		return endedErr(op.fn(), s.id)
	}
	return err
}

// do hands op to the handler goroutine and waits for its result. A cancelled
// task gives up; a write it was in the middle of ends the stream, whose client
// has part of it. cancel is nil for close, which a cancelled task must still be
// able to do.
func (s *streamState) do(op streamOp, cancel <-chan struct{}) error {
	op.done = make(chan error, 1)
	select {
	case s.ops <- op:
	case <-s.ended:
		return errStreamEnded
	case <-cancel:
		return runtime.ErrTaskCancelled()
	}
	select {
	case err := <-op.done:
		return err
	case <-cancel:
		s.cut("closed", "the task writing to it was cancelled")
		<-op.done
		return runtime.ErrTaskCancelled()
	}
}

// writeFn implements `httpd.write(stream, data)`: data (string or bytes) goes
// to the client as it is, buffered until flush, close or a few KiB.
func writeFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "httpd.write"
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 2 arguments (httpd.Stream, data), got %d", fn, len(args))
	}
	var data []byte
	switch args[1].Kind {
	case runtime.KindString:
		data = []byte(args[1].Str())
	case runtime.KindBytes:
		data = args[1].Bytes() // read only until do returns
	default:
		return runtime.Null(), fmt.Errorf("%s: data must be string or bytes, got %s", fn, args[1].Kind)
	}
	s, _, err := openStream(fn, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.Null(), s.send(streamOp{kind: opWrite, data: data}, ctx.Cancel.CancelSignal())
}

// flushFn implements `httpd.flush(stream)`: send what write has buffered.
func flushFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "httpd.flush"
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument (httpd.Stream), got %d", fn, len(args))
	}
	s, _, err := openStream(fn, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.Null(), s.send(streamOp{kind: opFlush}, ctx.Cancel.CancelSignal())
}

// closeFn implements `httpd.close(stream)`: flush and end the response. It
// throws when the response did not get out whole and no earlier call has said
// so; a second close does nothing.
func closeFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "httpd.close"
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument (httpd.Stream), got %d", fn, len(args))
	}
	id, err := extractID(fn, "Stream", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if id == 0 {
		return runtime.Null(), endedErr(fn, id)
	}
	streamsMu.Lock()
	s := streams[id]
	streamsMu.Unlock()
	if s != nil {
		if err := s.do(streamOp{kind: opClose}, nil); err != errStreamEnded {
			if err != nil && s.isCut() {
				tellEnded(id)
			}
			return runtime.Null(), err
		}
	}
	if end := tellEnded(id); end != nil {
		return runtime.Null(), end.err(fn)
	}
	return runtime.Null(), nil
}

// tellEnded returns why stream id ended if no call has said so yet. The record
// stays, for httpd.streamEnded.
func tellEnded(id int64) *streamEnd {
	streamsMu.Lock()
	defer streamsMu.Unlock()
	end := endedStreams[id]
	if end == nil || end.told {
		return nil
	}
	end.told = true
	return end
}

// streamEndedFn implements `httpd.streamEnded(stream) -> string`: the kind of
// the error that ended the stream ("closed", "timeout"), or "" while it is open
// and once the program closed it. A serve loop uses it to tell a client that
// left from an error of its handler.
func streamEndedFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "httpd.streamEnded"
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument (httpd.Stream), got %d", fn, len(args))
	}
	id, err := extractID(fn, "Stream", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	streamsMu.Lock()
	defer streamsMu.Unlock()
	if end := endedStreams[id]; end != nil {
		return runtime.StringVal(end.kind), nil
	}
	return runtime.StringVal(""), nil
}

// streamSetting reads the (httpd.Stream, ms) of the two settings; none reports
// 0 or the largest int, which both mean no limit.
func streamSetting(fnName string, args []Value) (s *streamState, d time.Duration, none bool, err error) {
	if len(args) != 2 {
		return nil, 0, false, fmt.Errorf("%s expects 2 arguments (httpd.Stream, ms), got %d", fnName, len(args))
	}
	ms, err := takeIntArg(fnName, args, 1, "ms")
	if err != nil {
		return nil, 0, false, err
	}
	if ms < 0 {
		return nil, 0, false, fmt.Errorf("%s: ms must be >= 0 (0 or %d = none), got %d", fnName, int64(math.MaxInt64), ms)
	}
	s, _, err = openStream(fnName, args[0])
	if err != nil {
		return nil, 0, false, err
	}
	if ms > int64(math.MaxInt64/time.Millisecond) {
		return s, 0, true, nil // about 292 years, or none
	}
	return s, time.Duration(ms) * time.Millisecond, ms == 0, nil
}

// setWriteDeadlineFn implements `httpd.setWriteDeadline(stream, ms)`: the whole
// stream ends ms from now, a blocked write included.
func setWriteDeadlineFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	s, d, none, err := streamSetting("httpd.setWriteDeadline", args)
	if err != nil {
		return runtime.Null(), err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deadline != nil {
		s.deadline.Stop()
		s.deadline = nil
	}
	if !none && !s.over {
		s.deadline = time.AfterFunc(d, func() { s.cut("timeout", "the write deadline passed") })
	}
	return runtime.Null(), nil
}

// setIdleTimeoutFn implements `httpd.setIdleTimeout(stream, ms)`: a write that
// makes no progress for ms fails and ends the stream.
func setIdleTimeoutFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	s, d, none, err := streamSetting("httpd.setIdleTimeout", args)
	if err != nil {
		return runtime.Null(), err
	}
	if none {
		d = 0
	}
	s.mu.Lock()
	s.idle = d
	s.mu.Unlock()
	return runtime.Null(), nil
}

// -------- upgrade --------

// upgradeState is a request for the handler goroutine to hand the connection
// over; result receives the outcome.
type upgradeState struct {
	status  int
	headers http.Header
	result  chan upgradeResult
}

type upgradeResult struct {
	conn Value
	err  error
}

// upgradeFn implements `httpd.upgrade(req, status, headers) -> net.Conn`: it
// sends the response head and hands the connection to the program.
func upgradeFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "httpd.upgrade"
	rs, status, headers, err := answerArgs(fn, args)
	if err != nil {
		return runtime.Null(), err
	}
	if !rs.r.ProtoAtLeast(1, 1) || rs.r.ProtoMajor != 1 {
		return runtime.Null(), fmt.Errorf("%s: only an HTTP/1.1 connection can be upgraded, this request came over %s", fn, rs.r.Proto)
	}
	rs.mu.Lock()
	all := append(append([]respHeader(nil), rs.respHeaders...), headers...)
	rs.mu.Unlock()
	head := http.Header{}
	applyHeaders(head, all)
	if _, ok := head["Content-Length"]; ok {
		return runtime.Null(), fmt.Errorf("%s: a %d response has no body, so no Content-Length", fn, status)
	}
	// The client reads what follows the head as the new protocol only when it
	// asked for that; to any other client it would be the next response.
	switch {
	case status == http.StatusSwitchingProtocols:
		proto := head.Get("Upgrade")
		if proto == "" {
			return runtime.Null(), fmt.Errorf("%s: a 101 response needs an Upgrade header naming the protocol", fn)
		}
		if !offered(rs.r.Header, proto) {
			return runtime.Null(), fmt.Errorf("%s: the request does not ask to upgrade to %q", fn, proto)
		}
		if !headerListHas(head.Values("Connection"), "upgrade") {
			head.Add("Connection", "Upgrade")
		}
	case status >= 200 && status <= 299 && rs.r.Method == http.MethodConnect:
	default:
		return runtime.Null(), fmt.Errorf("%s: status must be 101, or 200 to 299 for a CONNECT request, got %d for %s", fn, status, rs.r.Method)
	}
	u := &upgradeState{status: int(status), headers: head, result: make(chan upgradeResult, 1)}
	if err := rs.claim(fn, func() { rs.upgrade = u }); err != nil {
		return runtime.Null(), err
	}
	res := <-u.result // bounded by the head's write timeout
	return res.conn, res.err
}

// offered reports whether the request asks to upgrade to proto: every protocol
// proto names is in its Upgrade header, and Connection lists upgrade.
func offered(req http.Header, proto string) bool {
	if !headerListHas(req.Values("Connection"), "upgrade") {
		return false
	}
	for _, p := range strings.Split(proto, ",") {
		if !headerListHas(req.Values("Upgrade"), strings.TrimSpace(p)) {
			return false
		}
	}
	return true
}

// headerListHas reports whether a comma-separated header has the token,
// whatever its case.
func headerListHas(values []string, token string) bool {
	for _, v := range values {
		for _, p := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(p), token) {
				return true
			}
		}
	}
	return false
}

// serveUpgrade takes the connection from net/http, on the handler goroutine,
// and registers it with the net library. Its place under maxStreams is free
// again once the program closes it.
func (st *serverState) serveUpgrade(w http.ResponseWriter, rc *http.ResponseController, u *upgradeState) {
	const fn = "httpd.upgrade"
	c, buf, err := rc.Hijack()
	if err != nil {
		st.freeStream()
		http.Error(w, "cannot upgrade the connection", http.StatusInternalServerError)
		u.result <- upgradeResult{err: fmt.Errorf("%s: %v", fn, err)}
		return
	}
	// What the client sent ahead belongs to the new protocol.
	ahead, _ := buf.Reader.Peek(buf.Reader.Buffered())
	c = plainConn(c)
	conn, drop, err := netlib.AdoptConn(fn, c, append([]byte(nil), ahead...), st.freeStream)
	if err != nil {
		u.result <- upgradeResult{err: err}
		return
	}
	var head strings.Builder
	fmt.Fprintf(&head, "HTTP/1.1 %03d %s\r\n", u.status, http.StatusText(u.status))
	_ = u.headers.Write(&head)
	head.WriteString("\r\n")
	_ = c.SetWriteDeadline(time.Now().Add(st.writeTimeout))
	if _, err := c.Write([]byte(head.String())); err != nil {
		drop()
		end := streamEnd{kind: "closed", msg: "the client closed the connection"}
		if errors.Is(err, os.ErrDeadlineExceeded) {
			end = streamEnd{kind: "timeout", msg: "write timed out: the client stopped reading"}
		}
		u.result <- upgradeResult{err: end.err(fn)}
		return
	}
	_ = c.SetDeadline(time.Time{})
	u.result <- upgradeResult{conn: conn}
}
